package delegate

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestCodexMemorySummaryProbe(t *testing.T) {
	home := evalOrAbs(t.TempDir())
	dir := filepath.Join(home, ".codex", "memories")
	path := filepath.Join(dir, "memory_summary.md")
	policy := filepath.Join(t.TempDir(), "policy")
	check := func(status, want string) {
		t.Helper()
		recordMemoryProbe(policy, home, status)
		data, err := os.ReadFile(policy + ".probe")
		if err != nil {
			t.Fatal(err)
		}
		var p map[string]string
		if err = json.Unmarshal(data, &p); err != nil || len(p) != 3 || p["summary"] != want || p["runtime"] != status || strings.Contains(string(data), "private") || strings.Contains(string(data), home) {
			t.Fatal(string(data), err)
		}
		if _, err = time.Parse(time.RFC3339, p["checked_at"]); err != nil {
			t.Fatal(err)
		}
	}
	check("enabled", "absent")
	v2 := filepath.Join(home, ".codex", "memories_v2")
	if err := os.MkdirAll(v2, 0700); err != nil {
		t.Fatal(err)
	}
	v2Summary := filepath.Join(v2, "memory_summary.md")
	if err := os.WriteFile(v2Summary, []byte("private v2"), 0600); err != nil {
		t.Fatal(err)
	}
	check("enabled", "present")
	if err := os.Remove(v2Summary); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(policy+".probe", v2Summary); err != nil {
		t.Fatal(err)
	}
	check("enabled", "restricted")
	if err := os.Remove(v2Summary); err != nil {
		t.Fatal(err)
	}
	check("enabled", "absent")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	check("enabled", "absent")
	if err := os.WriteFile(path, []byte("private summary"), 0600); err != nil {
		t.Fatal(err)
	}
	check("enabled", "present")
	check("unsupported", "")
	if err := os.Rename(dir, dir+"-other"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir+"-other", dir); err != nil {
		t.Fatal(err)
	}
	check("enabled", "restricted")
}

func TestCodexMemoryGrantAndLaunch(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "seat-memory")
	home := filepath.Join(root, "session-homes", "secure", "codex-qa", "new")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, z := range []zone.Zone{zone.Secure, zone.Open} {
		if !slices.Contains(EffectiveDeniedReadPaths("", z, root, "", nil, nil), evalOrAbs(dir)) {
			t.Fatal("unprotected policy", z)
		}
	}
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	grant := filepath.Join(dir, fmt.Sprintf("grant-%x", sha256.Sum256([]byte(home))))
	key := strings.Repeat("b", 64)
	file := filepath.Join(dir, key)
	write(file, `{"native":true,"enabled":true}`)
	write(grant, "../outside")
	if memoryPolicy(root, home) != "" {
		t.Fatal("untrusted grant")
	}
	write(grant, key)
	if memoryPolicy(root, home) != file || memoryPolicy(root, home+"2") != "" {
		t.Fatal("incorrect scope")
	}
	write(grant+".owner", strings.Repeat("a", 64))
	if memoryPolicy(root, home) != "" {
		t.Fatal("different owner accepted")
	}
	write(grant+".owner", key)
	if memoryPolicy(root, home) != file {
		t.Fatal("owner not recognized")
	}
	write(file, `{"native":true,"enabled":false}`)
	if memoryPolicy(root, home) != "" {
		t.Fatal("disabled policy")
	}
	for _, argv := range [][]string{{"exec", "--sandbox", "read-only"}, (codexStrategy{}).residentArgs(nil, true)} {
		for _, probe := range []string{"", "memories unstable true", "external_agent_memory_import stable true", "memories stable false", "memories stable true"} {
			status := ""
			got := memoryFeatureArgs(probe, argv, &status)
			if status == "enabled" && !slices.Equal(got[:6], []string{"--enable", "memories", "-c", "features.external_agent_memory_import=false", "-c", "memories.dedicated_tools=true"}) {
				t.Fatal(got)
			}
			if !slices.Equal(got[len(got)-len(argv):], argv) || (status == "enabled") != (probe == "memories stable true") || (got[0] == "--enable") != (status == "enabled") {
				t.Fatal(got, status)
			}
			if status != "enabled" && got[1] != "features.memories=false" {
				t.Fatal(got)
			}
		}
	}
}
