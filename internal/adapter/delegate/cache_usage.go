package delegate

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sayaya1090/nerv/internal/port"
)

// Input accounting differs across providers. An absent counter is unknown, not zero.
func readCacheUsage(harness, raw string) *port.CacheUsage {
	var total *port.CacheUsage
	add := func(input, read int) {
		if read < 0 || input < read {
			return
		}
		if total == nil {
			total = &port.CacheUsage{}
		}
		total.InputTokens += input
		total.ReadTokens += read
	}
	scan := bufio.NewScanner(strings.NewReader(raw))
	scan.Buffer(make([]byte, 4096), maxDelegateCaptureBytes)
	for scan.Scan() {
		var e struct {
			Type  string
			Usage struct {
				Input    int  `json:"input_tokens"`
				Creation int  `json:"cache_creation_input_tokens"`
				Claude   *int `json:"cache_read_input_tokens"`
				Codex    *int `json:"cached_input_tokens"`
			}
			Data struct {
				Usage struct {
					In, Cached    int
					CacheReported bool
				}
			}
			Part struct {
				Tokens struct {
					Input int
					Cache struct {
						Read  *int
						Write int
					}
				}
			}
		}
		if json.Unmarshal(scan.Bytes(), &e) != nil {
			continue
		}
		u := e.Usage
		switch harness {
		case "claude":
			if e.Type == "result" && u.Claude != nil {
				add(u.Input+u.Creation+*u.Claude, *u.Claude)
			}

		case "codex":
			if e.Type == "turn.completed" && u.Codex != nil {
				add(u.Input, *u.Codex)
			}
		case "magi":
			v := e.Data.Usage
			if e.Type == "turn.finished" && v.CacheReported {
				add(v.In, v.Cached)
			}
		case "opencode":
			v := e.Part.Tokens
			if e.Type == "step_finish" && v.Cache.Read != nil {
				add(v.Input+v.Cache.Write+*v.Cache.Read, *v.Cache.Read)
			}
		}
	}
	return total
}

func agyTranscript(home, id string) string {
	if id == "" || id == "." || id == ".." || filepath.Base(id) != id {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity-cli", "brain", id, ".system_generated", "logs", "transcript.jsonl")
}

// The AGY stdout result includes input from previous turns. Its transcript reports
// uncached and cached tokens separately for each model step.
func agyTranscriptUsage(path string, offset int64) *port.CacheUsage {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if _, err = f.Seek(offset, io.SeekStart); err != nil {
		return nil
	}
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 4096), maxDelegateCaptureBytes)
	var result *port.CacheUsage
	seen := map[int]bool{}
	for scan.Scan() {
		var step struct {
			Index int  `json:"step_index"`
			Input *int `json:"input_tokens"`
			Read  *int `json:"cache_read_tokens"`
		}
		if json.Unmarshal(scan.Bytes(), &step) != nil || step.Input == nil || step.Read == nil || seen[step.Index] {
			continue
		}
		seen[step.Index] = true
		if result == nil {
			result = &port.CacheUsage{}
		}
		result.InputTokens += *step.Input + *step.Read
		result.ReadTokens += *step.Read
	}
	if scan.Err() != nil {
		return nil
	}
	return result
}
