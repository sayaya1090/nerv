package delegate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// The writable session home cannot grant itself access. A server-side grant
// belongs to one canonical session and must still point at an enabled policy.
func memoryPolicy(root, home string) string {
	if root == "" || home == "" {
		return ""
	}
	dir := filepath.Join(root, "seat-memory")
	if fi, e := os.Lstat(dir); e != nil || !fi.IsDir() {
		return ""
	}
	grant := filepath.Join(dir, fmt.Sprintf("grant-%x", sha256.Sum256([]byte(home))))
	if fi, err := os.Lstat(grant); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	b, err := os.ReadFile(grant)
	if err != nil || len(b) != 64 {
		return ""
	}
	if _, err = hex.DecodeString(string(b)); err != nil {
		return ""
	}
	// New grants bind the native store to the same workspace and seat
	// generation. Legacy grants have no owner until the next staged turn.
	if fi, err := os.Lstat(grant + ".owner"); !os.IsNotExist(err) {
		if err != nil || !fi.Mode().IsRegular() {
			return ""
		}
		if owner, err := os.ReadFile(grant + ".owner"); err != nil || string(owner) != string(b) {
			return ""
		}
	}
	file := filepath.Join(dir, string(b))
	if fi, err := os.Lstat(file); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	if _, err := os.Lstat(file + ".failed"); !os.IsNotExist(err) {
		return ""
	}
	data, err := os.ReadFile(file)
	var m struct{ Enabled, Native bool }
	if err != nil || json.Unmarshal(data, &m) != nil || !m.Enabled || !m.Native {
		return ""
	}
	return file
}

func codexMemoryFlags(ctx context.Context, bin string, spec SandboxSpec, env []string, dir string, policy string, args []string) []string {
	// Do not inherit an opt-in from a host config or enable on a failed probe.
	disabled := append([]string{"-c", "features.memories=false"}, args...)
	if policy == "" {
		return disabled
	}
	status := "restricted"
	defer func() { recordMemoryProbe(policy, spec.SandboxHome, status) }()
	// Check this exact binary under the same sandbox, including app-server
	// launches where the resident strategy replaces the original exec argv.
	wrapped, argv, err := WrapWithOSSandbox(bin, append(nativeMemoryArgs(), "features", "list"), spec)
	if err != nil {
		return disabled
	}
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probe, wrapped, argv...)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		if strings.Contains(string(out), "Unknown feature") {
			status = "unsupported"
		}
		return disabled
	}
	return memoryFeatureArgs(string(out), args, &status)
}

// Only record file presence at launch. A summary is not proof the model
// recalled it. Never follow a link or copy native memory into server state.
func codexSummaryState(home string) string {
	if home == "" || evalOrAbs(home) != home {
		return "restricted"
	}
	// Fresh profiles can use v2 while upgraded profiles retain v1.
	// Report file presence only, irrespective of which pipeline is active.
	state := "absent"
	for _, dir := range []string{"memories_v2", "memories"} {
		switch summaryFileState(home, dir) {
		case "restricted":
			return "restricted"
		case "present":
			state = "present"
		}
	}
	return state
}

func summaryFileState(home, dir string) string {
	path := home
	for _, part := range []string{".codex", dir, "memory_summary.md"} {
		path = filepath.Join(path, part)
		fi, err := os.Lstat(path)
		if os.IsNotExist(err) {
			return "absent"
		}
		if err != nil {
			return "restricted"
		}
		if part == "memory_summary.md" {
			if !fi.Mode().IsRegular() {
				return "restricted"
			}
			if fi.Size() > 0 {
				return "present"
			}
			return "absent"
		}
		if !fi.IsDir() {
			return "restricted"
		}
	}
	return "restricted"
}

func recordMemoryProbe(policy, home, status string) {
	summary := ""
	if status == "enabled" {
		summary = codexSummaryState(home)
	}
	data, _ := json.Marshal(map[string]string{"runtime": status, "summary": summary, "checked_at": time.Now().UTC().Format(time.RFC3339)})
	f, err := os.CreateTemp(filepath.Dir(policy), ".probe-*")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil && closeErr == nil {
		_ = os.Rename(f.Name(), policy+".probe")
	}
}

// Probe the same overrides used at launch. Dedicated tools allow scoped
// retrieval of individual summaries before global consolidation succeeds.
func nativeMemoryArgs() []string {
	return []string{"--enable", "memories", "-c", "features.external_agent_memory_import=false", "-c", "memories.dedicated_tools=true"}
}

func memoryFeatureArgs(output string, args []string, status *string) []string {
	*status = "unsupported"
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 3 && fields[0] == "memories" && fields[1] == "stable" && fields[2] == "true" {
			*status = "enabled"
			return append(nativeMemoryArgs(), args...)
		}
	}
	return append([]string{"-c", "features.memories=false"}, args...)
}
