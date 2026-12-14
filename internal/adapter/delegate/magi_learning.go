package delegate

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"regexp"
	"strings"
)

const routineStore = "dummy-plug.json"

var routinePartition = regexp.MustCompile(`^[a-f0-9]{64}\.json$`)

// The workspace session lock covers both startup and shutdown. Restrict all
// cleanup to real directories inside this home. Never follow a plugin link.
func scrubPluginStores(home string, keep bool) {
	root, err := os.OpenRoot(home)
	if err != nil {
		return
	}
	defer root.Close()
	for _, name := range []string{".magi-cfg", ".magi-data"} {
		base, err := statDir(root, name)
		if err != nil {
			continue
		}
		if !keep || !retainRoutineLearning(base) {
			_ = base.RemoveAll("plugin-data")
		}
		base.Close()
	}
}

func retainRoutineLearning(base *os.Root) bool {
	dir, err := statDir(base, "plugin-data")
	if err != nil {
		return false
	}
	defer dir.Close()
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return false
	}
	for _, e := range entries {
		switch e.Name() {
		case routineStore:
			if e.Type().IsRegular() && filterRoutineStore(dir) {
				continue
			}
		case routineStore + ".d":
			if e.IsDir() && retainRoutinePartitions(dir) {
				continue
			}
		}
		if dir.RemoveAll(e.Name()) != nil {
			return false
		}
	}
	return true
}

// Partitions contain the independently updated file, loop and code patterns.
// MAGI uses the SHA-256 of the observation key as the filename.
func retainRoutinePartitions(parent *os.Root) bool {
	dir, err := statDir(parent, routineStore+".d")
	if err != nil {
		return false
	}
	defer dir.Close()
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.Type().IsRegular() && routinePartition.MatchString(e.Name()) {
			continue
		}
		if dir.RemoveAll(e.Name()) != nil {
			return false
		}
	}
	return true
}

// Only learning keys survive. In particular, discard approvals, write
// receipts, generation delegations, scripts and provider settings.
func filterRoutineStore(dir *os.Root) bool {
	raw, err := dir.ReadFile(routineStore)
	var state map[string]json.RawMessage
	if err != nil || json.Unmarshal(raw, &state) != nil {
		return false
	}
	changed := false
	for k := range state {
		prefix, _, _ := strings.Cut(k, ":")
		switch prefix {
		case "routine_shapes", "routine_graph_index_v1", "routine_shell_dependencies",
			"routine_pipeline_families", "routine_inventory_edges_v2", "routine_loop",
			"routine_links_v2", "routine_saving", "routine_index", "routine_lifecycle",
			"routine_call_cost", "routine_code_terms", "routine_last_session":
			continue
		case "routine_trace":
			if cleanTrace(state[k]) {
				continue
			}
		case "routine_seen":
			// The next observation supplies the script again. Keep only its count.
			var seen map[string]struct {
				Count int `json:"count"`
			}
			if json.Unmarshal(state[k], &seen) == nil && len(seen) > 0 {
				cleaned, _ := json.Marshal(seen)
				changed = changed || !bytes.Equal(cleaned, state[k])
				state[k] = cleaned
				continue
			}
		case "routine_candidates":
			var candidates map[string]json.RawMessage
			if json.Unmarshal(state[k], &candidates) == nil {
				for id, c := range candidates {
					var meta struct{ Kind string }
					if json.Unmarshal(c, &meta) != nil || meta.Kind != "trace" || !cleanTrace(c) {
						delete(candidates, id)
						changed = true
					}
				}
				if len(candidates) > 0 {
					state[k], _ = json.Marshal(candidates)
					continue
				}
			}
		}
		delete(state, k)
		changed = true
	}
	if len(state) == 0 {
		return false
	}
	if !changed {
		return true
	}
	b, err := json.Marshal(state)
	if err != nil {
		return false
	}
	const tmp = ".nerv-learning.tmp"
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return false
	}
	defer dir.Remove(tmp)
	_, err = f.Write(b)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return false
	}
	return dir.Rename(tmp, routineStore) == nil
}

// Legacy traces kept prompts or raw arguments. Script candidates are excluded
// even if a record also claims to be an ordinary trace.
func cleanTrace(raw json.RawMessage) bool {
	var t struct {
		Prompt, Prompts, Script json.RawMessage
		Calls                   []struct{ Args json.RawMessage }
	}
	if json.Unmarshal(raw, &t) != nil || t.Prompt != nil || t.Prompts != nil || t.Script != nil {
		return false
	}
	for _, c := range t.Calls {
		if c.Args != nil {
			return false
		}
	}
	return true
}
