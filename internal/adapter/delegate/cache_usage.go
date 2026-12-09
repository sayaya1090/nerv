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
	var lastClaudeStepIn int
	var lastMagiStepIn int
	add := func(input, read, output, lastIn int) {
		if read < 0 || input < read {
			return
		}
		if total == nil {
			total = &port.CacheUsage{}
		}
		total.InputTokens += input
		total.ReadTokens += read
		if output > 0 {
			total.OutputTokens += output
		}
		if lastIn > 0 {
			total.LastInputTokens = lastIn
		}
	}
	scan := bufio.NewScanner(strings.NewReader(raw))
	scan.Buffer(make([]byte, 4096), maxDelegateCaptureBytes)
	for scan.Scan() {
		var e struct {
			Type    string
			Message struct {
				Usage struct {
					Input    int `json:"input_tokens"`
					Creation int `json:"cache_creation_input_tokens"`
					Read     int `json:"cache_read_input_tokens"`
				} `json:"usage"`
			} `json:"message"`
			Usage struct {
				Input    int  `json:"input_tokens"`
				Output   int  `json:"output_tokens"`
				Creation int  `json:"cache_creation_input_tokens"`
				Claude   *int `json:"cache_read_input_tokens"`
				Codex    *int `json:"cached_input_tokens"`
			}
			Data struct {
				Usage struct {
					In             int  `json:"in"`
					Out            int  `json:"out"`
					Cached         int  `json:"cached"`
					CacheReported  bool `json:"cacheReported"`
					LastIn         int  `json:"lastIn"`
					LastInSnake    int  `json:"last_in"`
					ContextTokens  int  `json:"contextTokens"`
					ContextTokensS int  `json:"context_tokens"`
				} `json:"usage"`
				ContextTokens  int `json:"contextTokens"`
				ContextTokensS int `json:"context_tokens"`
			} `json:"data"`
			Part struct {
				Tokens struct {
					Input  int
					Output int
					Cache  struct {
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
			if e.Type == "assistant" {
				mu := e.Message.Usage
				if stepIn := mu.Input + mu.Creation + mu.Read; stepIn > 0 {
					lastClaudeStepIn = stepIn
				}
			}
			if e.Type == "result" && u.Claude != nil {
				totIn := u.Input + u.Creation + *u.Claude
				lastIn := lastClaudeStepIn
				if lastIn == 0 {
					lastIn = totIn
				}
				add(totIn, *u.Claude, u.Output, lastIn)
			}

		case "codex":
			if e.Type == "turn.completed" && u.Codex != nil {
				add(u.Input, *u.Codex, u.Output, u.Input)
			}
		case "magi":
			v := e.Data.Usage
			explicitCtx := firstPositiveInt(v.LastIn, v.LastInSnake, v.ContextTokens, v.ContextTokensS, e.Data.ContextTokens, e.Data.ContextTokensS)
			switch e.Type {
			case "step.finished", "usage.updated", "turn.usage", "message.finished", "part.appended":
				stepIn := explicitCtx
				if stepIn == 0 {
					stepIn = v.In
				}
				if stepIn > 0 {
					lastMagiStepIn = stepIn
				}
			case "turn.finished":
				if v.CacheReported {
					lastIn := explicitCtx
					if lastIn == 0 {
						lastIn = lastMagiStepIn
					}
					if lastIn == 0 {
						lastIn = v.In
					}
					add(v.In, v.Cached, v.Out, lastIn)
				}
				lastMagiStepIn = 0
			}
		case "opencode":
			v := e.Part.Tokens
			if e.Type == "step_finish" && v.Cache.Read != nil {
				stepIn := v.Input + v.Cache.Write + *v.Cache.Read
				add(stepIn, *v.Cache.Read, v.Output, stepIn)
			}
		}
	}
	return total
}

func firstPositiveInt(vals ...int) int {
	for _, v := range vals {
		if v > 0 {
			return v
		}
	}
	return 0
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
			Index  int  `json:"step_index"`
			Input  *int `json:"input_tokens"`
			Read   *int `json:"cache_read_tokens"`
			Output *int `json:"output_tokens"`
		}
		if json.Unmarshal(scan.Bytes(), &step) != nil || step.Input == nil || step.Read == nil || seen[step.Index] {
			continue
		}
		seen[step.Index] = true
		if result == nil {
			result = &port.CacheUsage{}
		}
		stepIn := *step.Input + *step.Read
		result.InputTokens += stepIn
		result.ReadTokens += *step.Read
		if stepIn > 0 {
			result.LastInputTokens = stepIn
		}
		if step.Output != nil && *step.Output > 0 {
			result.OutputTokens += *step.Output
		}
	}
	if scan.Err() != nil {
		return nil
	}
	return result
}
