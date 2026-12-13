package delegate

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sayaya1090/nerv/internal/port"
)

type liveClaudeStepUsage struct {
	total, in, read, out int
}

// liveUsageTracker incrementally parses per-step token and cache usage from JSONL
// harness stdout streams (Magi, Claude, OpenCode, Codex) so NERV can report live
// context gauge updates via port.ReportLiveUsage during long turns.
type liveUsageTracker struct {
	harness           string
	magiSteps         port.CacheUsage
	magiAllCacheKnown bool
	claudeByMsg       map[string]liveClaudeStepUsage
	claudeSeq         int
	lastClaudeStepIn  int
	opencodeSteps     port.CacheUsage
	codexSteps        port.CacheUsage
}

func newLiveUsageTracker(harness string) *liveUsageTracker {
	return &liveUsageTracker{
		harness:           strings.ToLower(strings.TrimSpace(harness)),
		magiAllCacheKnown: true,
		claudeByMsg:       make(map[string]liveClaudeStepUsage),
	}
}

// LastClaudeInputTokens returns the last observed Claude per-step input token count
// (including cache creation + cache read) so resident post-turn normalization can preserve
// accurate context-window sizing.
func (t *liveUsageTracker) LastClaudeInputTokens() int {
	if t == nil {
		return 0
	}
	return t.lastClaudeStepIn
}

// FeedLine inspects one raw JSONL line from a harness stream and returns updated
// (totalTokens, cacheUsage, true) whenever step-level usage advances.
func (t *liveUsageTracker) FeedLine(rawLine string) (int, *port.CacheUsage, bool) {
	if t == nil {
		return 0, nil, false
	}
	trimmed := strings.TrimSpace(rawLine)
	if !strings.HasPrefix(trimmed, "{") || (!strings.Contains(trimmed, `"usage"`) && !strings.Contains(trimmed, `"tokens"`)) {
		return 0, nil, false
	}
	switch t.harness {
	case "magi":
		return t.feedMagi(trimmed)
	case "claude":
		return t.feedClaude(trimmed)
	case "opencode":
		return t.feedOpenCode(trimmed)
	case "codex":
		return t.feedCodex(trimmed)
	default:
		return 0, nil, false
	}
}

func (t *liveUsageTracker) feedMagi(line string) (int, *port.CacheUsage, bool) {
	var ev struct {
		Type string `json:"type"`
		Data struct {
			Usage struct {
				In            int  `json:"in"`
				Out           int  `json:"out"`
				Cached        int  `json:"cached"`
				CacheReported bool `json:"cacheReported"`
			} `json:"usage"`
		} `json:"data"`
	}
	if json.Unmarshal([]byte(line), &ev) != nil {
		return 0, nil, false
	}
	u := ev.Data.Usage
	switch ev.Type {
	case "step.finished":
		if u.In <= 0 && u.Out <= 0 {
			return 0, nil, false
		}
		t.magiSteps.InputTokens += u.In
		t.magiSteps.OutputTokens += u.Out
		t.magiSteps.ReadTokens += u.Cached
		if u.In > 0 {
			t.magiSteps.LastInputTokens = u.In
		}
		t.magiAllCacheKnown = t.magiAllCacheKnown && (u.CacheReported || u.Cached > 0)
		var cache *port.CacheUsage
		if t.magiAllCacheKnown {
			cp := t.magiSteps
			cache = &cp
		}
		return t.magiSteps.InputTokens + t.magiSteps.OutputTokens, cache, true
	case "usage.updated", "turn.usage", "turn.finished":
		tot := u.In + u.Out
		if tot <= 0 {
			return 0, nil, false
		}
		var cache *port.CacheUsage
		if u.CacheReported || u.Cached > 0 {
			cache = &port.CacheUsage{
				InputTokens:     u.In,
				OutputTokens:    u.Out,
				ReadTokens:      u.Cached,
				LastInputTokens: firstPositiveInt(t.magiSteps.LastInputTokens, u.In),
			}
		}
		return tot, cache, true
	default:
		return 0, nil, false
	}
}

func (t *liveUsageTracker) feedClaude(line string) (int, *port.CacheUsage, bool) {
	var ev struct {
		Type    string `json:"type"`
		Message struct {
			ID    string `json:"id"`
			Usage struct {
				InputTokens              int `json:"input_tokens"`
				CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
				CacheReadInputTokens     int `json:"cache_read_input_tokens"`
				OutputTokens             int `json:"output_tokens"`
			} `json:"usage"`
		} `json:"message"`
		Usage struct {
			InputTokens              int `json:"input_tokens"`
			CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
			CacheReadInputTokens     int `json:"cache_read_input_tokens"`
			OutputTokens             int `json:"output_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal([]byte(line), &ev) != nil {
		return 0, nil, false
	}
	switch ev.Type {
	case "assistant":
		u := ev.Message.Usage
		stepIn := u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
		tot := stepIn + u.OutputTokens
		if tot <= 0 {
			return 0, nil, false
		}
		key := ev.Message.ID
		if key == "" {
			t.claudeSeq++
			key = fmt.Sprintf("anon-%d", t.claudeSeq)
		}
		t.claudeByMsg[key] = liveClaudeStepUsage{
			total: tot,
			in:    stepIn,
			read:  u.CacheReadInputTokens,
			out:   u.OutputTokens,
		}
		if stepIn > 0 {
			t.lastClaudeStepIn = stepIn
		}
		var sumTot, sumIn, sumRead, sumOut int
		for _, s := range t.claudeByMsg {
			sumTot += s.total
			sumIn += s.in
			sumRead += s.read
			sumOut += s.out
		}
		var cu *port.CacheUsage
		if sumIn > 0 {
			cu = &port.CacheUsage{
				InputTokens:     sumIn,
				ReadTokens:      sumRead,
				OutputTokens:    sumOut,
				LastInputTokens: t.lastClaudeStepIn,
			}
		}
		return sumTot, cu, true
	case "result":
		u := ev.Usage
		in := u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
		tot := in + u.OutputTokens
		if tot <= 0 {
			return 0, nil, false
		}
		var cu *port.CacheUsage
		if in > 0 {
			cu = &port.CacheUsage{
				InputTokens:     in,
				ReadTokens:      u.CacheReadInputTokens,
				OutputTokens:    u.OutputTokens,
				LastInputTokens: firstPositiveInt(t.lastClaudeStepIn, in),
			}
		}
		return tot, cu, true
	default:
		return 0, nil, false
	}
}

func (t *liveUsageTracker) feedOpenCode(line string) (int, *port.CacheUsage, bool) {
	var ev struct {
		Type string `json:"type"`
		Part struct {
			Tokens struct {
				Input  int `json:"input"`
				Output int `json:"output"`
				Cache  struct {
					Read  int `json:"read"`
					Write int `json:"write"`
				} `json:"cache"`
			} `json:"tokens"`
		} `json:"part"`
	}
	if json.Unmarshal([]byte(line), &ev) != nil {
		return 0, nil, false
	}
	tk := ev.Part.Tokens
	stepIn := tk.Input + tk.Cache.Read + tk.Cache.Write
	if stepIn <= 0 && tk.Output <= 0 {
		return 0, nil, false
	}
	t.opencodeSteps.InputTokens += stepIn
	t.opencodeSteps.ReadTokens += tk.Cache.Read
	t.opencodeSteps.OutputTokens += tk.Output
	if stepIn > 0 {
		t.opencodeSteps.LastInputTokens = stepIn
	}
	cp := t.opencodeSteps
	return cp.InputTokens + cp.OutputTokens, &cp, true
}

func (t *liveUsageTracker) feedCodex(line string) (int, *port.CacheUsage, bool) {
	var ev struct {
		Type  string `json:"type"`
		Usage struct {
			InputTokens       int `json:"input_tokens"`
			CachedInputTokens int `json:"cached_input_tokens"`
			OutputTokens      int `json:"output_tokens"`
			TotalTokens       int `json:"total_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal([]byte(line), &ev) != nil {
		return 0, nil, false
	}
	u := ev.Usage
	if u.InputTokens <= 0 && u.OutputTokens <= 0 && u.TotalTokens <= 0 {
		return 0, nil, false
	}
	t.codexSteps.InputTokens += u.InputTokens
	t.codexSteps.ReadTokens += u.CachedInputTokens
	outTok := u.OutputTokens
	if outTok == 0 && u.TotalTokens > u.InputTokens {
		outTok = u.TotalTokens - u.InputTokens
	}
	t.codexSteps.OutputTokens += outTok
	if u.InputTokens > 0 {
		t.codexSteps.LastInputTokens = u.InputTokens
	}
	cp := t.codexSteps
	return cp.InputTokens + cp.OutputTokens, &cp, true
}
